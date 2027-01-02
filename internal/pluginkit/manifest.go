// Package pluginkit defines WeManageIt plugins: the manifest a plugin ships,
// how it is checked, packed into a bundle, and listed in a signed catalog.
// It has no server dependencies, so Core and the wmi CLI share it.
package pluginkit

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// API is the newest plugin API version this Core implements. Older
// versions are still accepted: version 2 adds permissions (WeManageIt
// operations), agent fields and egress through an agent; version 3 adds
// what lets a plugin extend Core (see contributes.go); version 4 adds
// charts, row details, events, Flow steps and files (see api4.go);
// version 5 adds richer fields and results, paged tables and capabilities
// (see api5.go); version 6 adds workspaces, scopes, approvals, Core-held
// credentials and contributions to Core's own features (see api6.go);
// version 7 adds Builder nodes, credential types and icons (see api7.go);
// version 8 adds Notifications event types, sources, providers and
// templates (see api8.go); version 9 adds the workspace area a plugin's
// page suggests appearing in (see area.go); version 10 adds a path to
// Core-held credentials and a switch that lets a typed address be private
// (see api10.go); version 11 adds guarded actions: plugin rights, a switch
// per action, the Change Calendar, audited inputs and capped lists (see
// api11.go).
// API 13 adds a panel on Work issues (contributes.workIssuePanel).
// API 14 adds publishing through a reverse proxy and mesh evidence for
// Network Paths (contributes.publish and contributes.mesh, see api14.go).
// API 15 adds 32 rights, console ports set per connection and connection
// fields guarded like the actions they steer, the caller's email for a
// guarded action that asks, and inputs an approval hides (see api15.go).
// API 16 adds Work field types, card badges, gadgets and request forms (see
// api16.go).
// API 17 adds Flow templates a plugin ships, backup state a plugin reads,
// a form-login credential type and wider tables searched per connection
// (see api17.go).
// API 18 lets an event type be a change in WeManageIt's change timeline
// (events[].change, see api18.go).
// API 20 adds folders a connection names on a server (folders.go) and
// tools the assistant, MCP clients and the CLI may run (tools.go). 19 was never released.
// API 21 adds a tour of the plugin's page (tour.go).
// API 22 adds DHCP leases and DNS records for the network inventory (see
// network.go).
// API 23 adds ways to rotate a provider's token for Secrets Management
// (see api23.go).
// API 24 adds registering apps with an identity provider (see signon.go)
// and the backup state of the containers that run a plugin's own apps
// (ctx.backups.apps, with host backups.read and contributes.apps), and
// tenancy, how tenants use the plugin (tenancy24.go).
// API 25 adds a workspace area of the plugin's own and sections that show a
// page of the connected service in a frame (api25.go).
// API 28 adds a panel on a person's page under Identity & Access (api28.go).
const API = 28

// ManifestFile is the manifest's name at the root of a plugin.
const ManifestFile = "plugin.json"

// Manifest describes a plugin: who made it, what it connects to, the
// Integrations page it adds and the handlers that page calls.
type Manifest struct {
	// Schema is the JSON Schema editors check plugin.json against
	// (plugin.schema.json); Core ignores it.
	Schema      string `json:"$schema,omitempty"`
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Publisher   string `json:"publisher"`
	Summary     string `json:"summary"`
	Description string `json:"description,omitempty"`
	Category    string `json:"category"`
	License     string `json:"license"`
	Homepage    string `json:"homepage,omitempty"`
	// API is the plugin API version the plugin was written for.
	API        int        `json:"api"`
	Connection Connection `json:"connection"`
	// Egress lists the only hosts handlers may reach: a host or host:port,
	// or {field} for the host of a url field in the connection. Either may
	// end in "via {field}", naming an agent field: when the administrator
	// chooses a server there, requests to the host are relayed through that
	// server's agent (API 2).
	Egress []string `json:"egress"`
	// Permissions are what the plugin may do in WeManageIt itself (API 2).
	Permissions *Permissions       `json:"permissions,omitempty"`
	Page        *Page              `json:"page,omitempty"`
	Handlers    map[string]Handler `json:"handlers"`
	// Host, Schedules, Startup, Hooks and Contributes extend Core (API 3).
	Host      []string   `json:"host,omitempty"`
	Schedules []Schedule `json:"schedules,omitempty"`
	Startup   string     `json:"startup,omitempty"`
	// Install runs once after the plugin is installed or updated, before it
	// has a connection, as part of the install's Execution.
	Install     string       `json:"install,omitempty"`
	Hooks       []Hook       `json:"hooks,omitempty"`
	Contributes *Contributes `json:"contributes,omitempty"`
	// Events are what the plugin reports happening in its service, and
	// Sources where Core gets them: a polling handler or a webhook Core
	// authenticates (API 4).
	Events  []Event  `json:"events,omitempty"`
	Sources []Source `json:"sources,omitempty"`
	// Icon, Credentials and Nodes add the plugin to the Flow Builder: its
	// icon (an .svg in the bundle or lucide:<name>), credential types and
	// nodes (API 7).
	Icon        string           `json:"icon,omitempty"`
	Credentials []CredentialType `json:"credentials,omitempty"`
	Nodes       []Node           `json:"nodes,omitempty"`
	// Area is the workspace area the plugin suggests its page appears in
	// besides Integrations, by id (Areas); an administrator may choose
	// another (API 9, area.go).
	Area string `json:"area,omitempty"`
	// OwnArea makes the page a workspace area of its own, with area "own"
	// (API 25, api25.go).
	OwnArea *OwnArea `json:"ownArea,omitempty"`
	// Keywords are other words people search the Marketplace for, such as
	// "ssl" for a certificate service (API 9, categories.go).
	Keywords []string `json:"keywords,omitempty"`
	// Rights are the plugin's own rights, which its handlers may require
	// (API 11, api11.go).
	Rights []PluginRight `json:"rights,omitempty"`
	// Consoles are live consoles Core relays to the browser (API 12,
	// api12.go).
	Consoles []Console `json:"consoles,omitempty"`
	// Tenancy says how tenants use the plugin; none is platform only (API
	// 24, tenancy24.go).
	Tenancy *Tenancy `json:"tenancy,omitempty"`
	// code is the bundle's SHA-256: the manifest's own digest does not
	// change with the handlers.
	code string
}

// Code is the SHA-256 of the bundle the manifest came in, empty when it
// came in none.
func (m *Manifest) Code() string { return m.code }

// From notes it for a manifest that was stored apart from its bundle.
func (m *Manifest) From(sha256 string) { m.code = sha256 }

// Permissions name the WeManageIt API operations handlers may call, by the
// names wmi ops lists. Each call acts as the administrator using the plugin
// and is limited to these operations.
type Permissions struct {
	Operations []string `json:"operations,omitempty"`
}

// Route is where a handler's request to a host goes: straight out, or
// through the agent of the environment Via names.
type Route struct {
	Host string
	Via  string
	// Pin is the SHA-256 fingerprint of the only certificate trusted for
	// the host (API 4); Core makes the requests.
	Pin string
}

// Connection is the setup panel: the fields an administrator fills in, and
// the read handler that tests them.
type Connection struct {
	Fields []Field `json:"fields"`
	Test   string  `json:"test,omitempty"`
	// Multiple allows several named connections (API 3).
	Multiple bool `json:"multiple,omitempty"`
	// Scopes split a connection into parts bound to workspaces, and Auth
	// are credentials Core holds and adds on egress (API 6, api6.go).
	Scopes *Scopes `json:"scopes,omitempty"`
	Auth   []Auth  `json:"auth,omitempty"`
	// Share offers fields to Core data sources of one kind (API 6).
	Share *Share `json:"share,omitempty"`
	// Folders are folders or files on a server that handlers may use
	// through ctx.files (API 20, folders.go).
	Folders []Folder `json:"folders,omitempty"`
}

// Field is one input: in the setup panel, or asked for by an action.
type Field struct {
	ID          string   `json:"id"`
	Label       string   `json:"label"`
	Type        string   `json:"type"`
	Required    bool     `json:"required,omitempty"`
	Hint        string   `json:"hint,omitempty"`
	Placeholder string   `json:"placeholder,omitempty"`
	Options     []Option `json:"options,omitempty"`
	Default     any      `json:"default,omitempty"`
	// OptionsFrom is a read handler returning a select's options as
	// [{value, label}], for choices only the service knows (API 3).
	OptionsFrom string `json:"optionsFrom,omitempty"`
	// API 5 (see api5.go): a select taking several values, its options
	// searched by the optionsFrom handler, and fixed input for it; when
	// the field shows; a list's item fields and bounds; a code field's
	// language; a file field's accepted types and size.
	Multiple    bool             `json:"multiple,omitempty"`
	Search      bool             `json:"search,omitempty"`
	OptionsArgs map[string]any   `json:"optionsArgs,omitempty"`
	When        map[string]Match `json:"when,omitempty"`
	Fields      []Field          `json:"fields,omitempty"`
	Min         int              `json:"min,omitempty"`
	Max         int              `json:"max,omitempty"`
	Language    string           `json:"language,omitempty"`
	Accept      string           `json:"accept,omitempty"`
	MaxBytes    int              `json:"maxBytes,omitempty"`
	// AllowAll lets a cidr field take 0.0.0.0/0 and ::/0 (API 6).
	AllowAll bool `json:"allowAll,omitempty"`
	// Private names a boolean connection field: this url field's address
	// may be on a private network only while that field is on (API 10,
	// api10.go). Without it, an address an administrator typed may be.
	Private string `json:"private,omitempty"`
	// Guards names handlers whose guards a change to this connection field
	// needs, because the field decides what those handlers do (API 15,
	// api15.go).
	Guards []string `json:"guards,omitempty"`
	// Confirms marks an action's or form's text field as a typed
	// confirmation, such as the email of the user an action changes: only
	// such a field may be among the inputs an approval hides (API 15).
	Confirms bool `json:"confirms,omitempty"`
}

// Option is one choice of a select field.
type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// Handler is an exported function in one of the plugin's files. Read
// handlers fill views; write handlers change things and are recorded.
type Handler struct {
	File   string `json:"file"`
	Export string `json:"export"`
	Mode   string `json:"mode"`
	Label  string `json:"label,omitempty"`
	// Timeout bounds a job handler, in seconds; StepUp requires a recent
	// sign-in before the handler runs (API 3).
	Timeout int  `json:"timeout,omitempty"`
	StepUp  bool `json:"stepUp,omitempty"`
	// Approval makes a call wait for someone else's approval, and
	// WorkspaceRole is the least workspace role that may call it on a
	// workspace's connection (API 6).
	Approval      *Approval `json:"approval,omitempty"`
	WorkspaceRole string    `json:"workspaceRole,omitempty"`
	// TenantRole opens the handler to the tenants the plugin is on for:
	// the least role there that may call it (API 24, tenancy24.go).
	TenantRole string `json:"tenantRole,omitempty"`
	// Right, EnabledBy, Change, Audit and Bulk guard an action Core runs:
	// a right the caller must hold, a boolean connection field that must
	// be on, a Change Calendar check, inputs recorded in the audit trail,
	// and a cap on an input list (API 11, api11.go).
	Right     string   `json:"right,omitempty"`
	EnabledBy string   `json:"enabledBy,omitempty"`
	Change    bool     `json:"change,omitempty"`
	Audit     []string `json:"audit,omitempty"`
	Bulk      *Bulk    `json:"bulk,omitempty"`
	// CallerEmail gives a guarded write handler the email address of the
	// person calling it, such as for a test email sent only to them (API
	// 15, api15.go). Installing or updating to it asks for consent.
	CallerEmail bool `json:"callerEmail,omitempty"`
}

// Page is the plugin's page under Integrations.
type Page struct {
	Title string `json:"title"`
	Tabs  []Tab  `json:"tabs"`
	// Capabilities is a read handler returning {flag: boolean} for the
	// connection, which tabs and sections may require (API 5).
	Capabilities string `json:"capabilities,omitempty"`
	// Tour is a short tour of the page (API 21, tour.go).
	Tour *Tour `json:"tour,omitempty"`
}

// Tab is one tab of the page, made of sections drawn by Core.
type Tab struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Sections []View `json:"sections"`
	// Icon is lucide:<name>, shown beside the tab in the sidebar of the
	// plugin's own area (API 25).
	Icon string `json:"icon,omitempty"`
	// Requires names a capability flag, or !flag, the tab needs (API 5).
	Requires string `json:"requires,omitempty"`
	// TenantsOnly leaves the tab out of the platform's page (API 24).
	TenantsOnly bool `json:"tenantsOnly,omitempty"`
	// Connections `all` shows a table's rows from every connection of a
	// plugin with several, with a Connection column; row actions and
	// details use the row's connection (API 17).
	Connections string `json:"connections,omitempty"`
}

// View is a section Core draws: a table or facts filled by a read handler,
// or a form that submits to a write handler.
type View struct {
	Type  string `json:"type"`
	Title string `json:"title,omitempty"`
	// Source is the read handler for a table or facts, and Args its input.
	Source string         `json:"source,omitempty"`
	Args   map[string]any `json:"args,omitempty"`
	// Filters are inputs above a table whose values join Args.
	Filters []Field `json:"filters,omitempty"`
	// Table: its columns, the field naming a row, whether it is searchable,
	// and actions on the whole table (Toolbar) or on a row (Actions).
	Columns []Column   `json:"columns,omitempty"`
	Key     string     `json:"key,omitempty"`
	Search  SearchMode `json:"search,omitempty"`
	Toolbar []Action   `json:"toolbar,omitempty"`
	Actions []Action   `json:"actions,omitempty"`
	Empty   string     `json:"empty,omitempty"`
	// Facts: the values shown.
	Items []Column `json:"items,omitempty"`
	// Form: its fields, the handler it submits to and its button. A read
	// handler's result is shown as text, such as an export.
	Fields  []Field `json:"fields,omitempty"`
	Handler string  `json:"handler,omitempty"`
	Submit  string  `json:"submit,omitempty"`
	Help    string  `json:"help,omitempty"`
	// Chart: line (time series) or bar, the row key on the x axis, one or
	// two series and the unit of their values (API 4).
	Chart  string   `json:"chart,omitempty"`
	X      string   `json:"x,omitempty"`
	Series []Series `json:"series,omitempty"`
	Unit   string   `json:"unit,omitempty"`
	// Detail opens one row of a table in a drawer drawn from sections
	// bound to the row (API 4).
	Detail *Detail `json:"detail,omitempty"`
	// Console names a declared console a console section shows (API 12).
	Console string `json:"console,omitempty"`
	// Address names the connection's url field whose pages a frame section
	// shows (API 25). Source answers which one.
	Address string `json:"address,omitempty"`
	// API 5: a table paged by its source; a form's starting values from a
	// read handler, and its danger and confirm; the capability flag, or
	// !flag, a section needs.
	Paging   string `json:"paging,omitempty"`
	PageSize int    `json:"pageSize,omitempty"`
	Values   string `json:"values,omitempty"`
	Danger   bool   `json:"danger,omitempty"`
	Confirm  string `json:"confirm,omitempty"`
	Requires string `json:"requires,omitempty"`
	// Connections `all` shows a table's rows from every connection of a
	// plugin with several, with a Connection column; row actions and
	// details use the row's connection (API 17).
	Connections string `json:"connections,omitempty"`
	// ConfirmText is what a form asks the person to type, such as
	// "{name}" (API 6).
	ConfirmText string `json:"confirmText,omitempty"`
	// API 24 (layout24.go): a table's rows as cards; how often, in seconds,
	// an open table or facts read again; the tab of a detail page the
	// section is on.
	Card    *Card  `json:"card,omitempty"`
	Refresh int    `json:"refresh,omitempty"`
	Tab     string `json:"tab,omitempty"`
}

// Column is a value in a table row or a fact. Tones colour a status: value
// to good, warn, bad or neutral; the words always show.
type Column struct {
	Key    string            `json:"key"`
	Label  string            `json:"label"`
	Format string            `json:"format,omitempty"`
	Tones  map[string]string `json:"tones,omitempty"`
}

// Action calls a write handler. Its input is Args, then the row values
// Bind names (input field to row key), then the Fields it asks for. When
// shows a row action only on rows whose values match (row key to value).
type Action struct {
	Label   string            `json:"label"`
	Handler string            `json:"handler"`
	Fields  []Field           `json:"fields,omitempty"`
	Args    map[string]any    `json:"args,omitempty"`
	Bind    map[string]string `json:"bind,omitempty"`
	When    map[string]string `json:"when,omitempty"`
	Confirm string            `json:"confirm,omitempty"`
	Danger  bool              `json:"danger,omitempty"`
	// API 5: Values starts a row action's fields at row values (field to
	// row key), and Then is what follows: refresh, open, replace or none.
	Values map[string]string `json:"values,omitempty"`
	Then   string            `json:"then,omitempty"`
	// ConfirmText is what the person types before a danger action runs,
	// such as "{name}" for the bound name (API 6).
	ConfirmText string `json:"confirmText,omitempty"`
}

var (
	idPattern      = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$`)
	versionPattern = regexp.MustCompile(`^(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})$`)
	namePattern    = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,63}$`)
	tabPattern     = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	// operationPattern matches the API operation names wmi ops lists.
	operationPattern = regexp.MustCompile(`^[a-z][A-Za-z0-9]{0,79}$`)
	hostPattern      = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)*(:[0-9]{1,5})?$`)
)

var fieldTypes = map[string]bool{"text": true, "url": true, "secret": true, "number": true, "select": true, "textarea": true, "boolean": true, "email": true}
var formats = map[string]bool{"": true, "text": true, "mono": true, "number": true, "bytes": true, "date": true, "status": true, "bool": true, "list": true, "link": true, "meter": true}
var tones = map[string]bool{"good": true, "warn": true, "bad": true, "neutral": true}

// Problems lists what is wrong with a manifest. files are the plugin's
// file names, so handlers must name a file it ships; nil skips that check.
func (m *Manifest) Problems(files map[string]bool) []string {
	var out []string
	bad := func(format string, a ...any) { out = append(out, fmt.Sprintf(format, a...)) }
	if len(m.ID) < 3 || len(m.ID) > 64 || !idPattern.MatchString(m.ID) {
		bad("id must be 3-64 lowercase letters, digits, dots and hyphens, such as dev.example.mailcow")
	}
	if !versionPattern.MatchString(m.Version) {
		bad("version must be major.minor.patch, such as 1.0.0")
	}
	text := func(name, v string, max int) {
		if strings.TrimSpace(v) == "" || len(v) > max {
			bad("%s is required, up to %d characters", name, max)
		}
	}
	text("name", m.Name, 60)
	text("publisher", m.Publisher, 80)
	text("summary", m.Summary, 160)
	text("license", m.License, 60)
	if len(m.Description) > 2000 {
		bad("description is up to 2000 characters")
	}
	// A category this Core does not know (a newer Core's) is shelved as
	// other rather than refused (categories.go).
	if !categoryPattern.MatchString(m.Category) {
		bad("category must be a lowercase id such as %s", strings.Join(Categories, ", "))
	} else if need := newCategories[m.Category]; m.API < need {
		bad("category %s needs api %d", m.Category, need)
	}
	m.keywordProblems(bad)
	if m.API < 1 || m.API > API {
		bad("api must be 1-%d; this WeManageIt implements plugin API %d", API, API)
	}
	if m.Permissions != nil {
		if m.API < 2 {
			bad("permissions need api 2")
		}
		if len(m.Permissions.Operations) > 100 {
			bad("permissions: up to 100 operations")
		}
		seen := map[string]bool{}
		for _, op := range m.Permissions.Operations {
			if !operationPattern.MatchString(op) || seen[op] {
				bad("permissions: operation %q must be a unique name as wmi ops lists it, such as listEnvironments", op)
			}
			seen[op] = true
		}
	}
	// An API 7 plugin of declarative nodes needs no code at all.
	if (len(m.Handlers) == 0 && !(m.API >= 7 && len(m.Nodes) > 0)) || len(m.Handlers) > 200 {
		bad("handlers: declare 1-200 handlers")
	}
	for name, h := range m.Handlers {
		if !namePattern.MatchString(name) {
			bad("handler %q: names start with a letter and use letters, digits and _", name)
		}
		if !validFile(h.File) {
			bad("handler %q: file must be a relative .ts or .js path inside the plugin", name)
		} else if files != nil && !files[h.File] {
			bad("handler %q: %s is not in the plugin", name, h.File)
		}
		if !namePattern.MatchString(h.Export) {
			bad("handler %q: export must name a function", name)
		}
		if h.Mode != "read" && h.Mode != "write" && h.Mode != "job" && h.Mode != "node" {
			bad("handler %q: mode must be read, write, job or node", name)
		}
	}
	handler := func(where, name, mode string) {
		h, ok := m.Handlers[name]
		switch {
		case !ok:
			bad("%s: handler %q is not declared", where, name)
		case mode == "write" && h.Mode == "job":
			// A job changes things too, as an Execution.
		case mode != "" && h.Mode != mode:
			bad("%s: handler %q must be a %s handler", where, name, mode)
		}
	}
	var fields func(where string, list []Field) map[string]Field
	fields = func(where string, list []Field) map[string]Field {
		seen := map[string]Field{}
		for _, f := range list {
			w := where + " field " + strconv.Quote(f.ID)
			if !namePattern.MatchString(f.ID) {
				bad("%s: ids start with a letter and use letters, digits and _", w)
			}
			if _, dup := seen[f.ID]; dup {
				bad("%s: duplicate id", w)
			}
			seen[f.ID] = f
			if strings.TrimSpace(f.Label) == "" {
				bad("%s: label is required", w)
			}
			switch {
			case f.Type == "agent" && where != "connection":
				bad("%s: agent fields belong in the connection", w)
			case f.Type == "agent" && m.API < 2:
				bad("%s: agent fields need api 2", w)
			case f.Type == "fingerprint" && (where != "connection" || m.API < 4):
				bad("%s: fingerprint fields belong in the connection, with api 4", w)
			case fieldTypes5[f.Type]:
				// Checked with the rest of API 5 below.
			case fieldTypes6[f.Type]:
				if m.API < 6 || where == "connection" {
					bad("%s: cidr fields need api 6, and belong in dialogs, forms, filters and Flow step inputs", w)
				}
			case !fieldTypes[f.Type] && f.Type != "agent" && f.Type != "fingerprint" && !(where == "connection" && connectionFieldTypes[f.Type]):
				bad("%s: type must be text, url, secret, number, select, textarea, boolean, email, list, code, file, cidr or agent", w)
			}
			if f.AllowAll && f.Type != "cidr" {
				bad("%s: allowAll is for cidr fields", w)
			}
			if f.Private != "" && (where != "connection" || f.Type != "url") {
				bad("%s: private is for url fields of the connection", w)
			}
			m.fieldProblems5(where, w, f, seen, handler, fields, bad)
			if f.OptionsFrom != "" {
				handler(w+" optionsFrom", f.OptionsFrom, "read")
				if f.Type != "select" || m.API < 3 {
					bad("%s: optionsFrom is for select fields, with api 3", w)
				}
			}
			if f.Type == "select" && len(f.Options) == 0 && f.OptionsFrom == "" {
				bad("%s: a select needs options", w)
			}
		}
		return seen
	}
	conn := fields("connection", m.Connection.Fields)
	if m.Connection.Test != "" {
		handler("connection test", m.Connection.Test, "read")
	}
	if len(m.Egress) > 20 {
		bad("egress: up to 20 hosts")
	}
	targets := map[string]bool{}
	for _, e := range m.Egress {
		if m.egress6(e, conn, targets, bad) {
			// API 6: a list's items, or a pattern of bounded values.
			continue
		}
		target, via, relayed := strings.Cut(e, " via ")
		if t, pin, pinned := strings.Cut(target, " pin "); pinned {
			// API 4: Core makes the requests, trusting only the
			// certificate whose fingerprint the field holds. With via
			// too ("{url} pin {fp} via {server}"), a connection sets one
			// of the two.
			target = t
			f, ok := conn[strings.Trim(pin, "{}")]
			switch {
			case m.API < 4:
				bad("egress %q: pin needs api 4", e)
			case !strings.HasPrefix(pin, "{") || !strings.HasSuffix(pin, "}") || !ok || f.Type != "fingerprint":
				bad("egress %q: pin {field} must name a fingerprint field of the connection, before any via", e)
			}
		}
		// One entry per host, so its route is never ambiguous.
		if targets[target] {
			bad("egress %q: %s is declared twice; combine its pin and via in one entry", e, target)
		}
		targets[target] = true
		if relayed {
			f, ok := conn[strings.Trim(via, "{}")]
			switch {
			case m.API < 2:
				bad("egress %q: via needs api 2", e)
			case !strings.HasPrefix(via, "{") || !strings.HasSuffix(via, "}") || !ok || f.Type != "agent":
				bad("egress %q: via {field} must name an agent field of the connection", e)
			}
		}
		if strings.HasPrefix(target, "*.") {
			// API 7: every host under a domain, for the requests Core
			// sends (declarative nodes and credential types), never a
			// handler's own.
			switch {
			case m.API < 7:
				bad("egress %q: *.domain needs api 7", e)
			case e != target:
				bad("egress %q: *.domain takes no pin or via", e)
			case !WildcardHost(target):
				bad("egress %q: *.domain names a domain under a top-level domain, such as *.amazonaws.com, without a port", e)
			}
		} else if strings.HasPrefix(target, "{") {
			f, ok := conn[strings.Trim(target, "{}")]
			if !strings.HasSuffix(target, "}") || !ok || f.Type != "url" {
				bad("egress %q: {field} must name a url field of the connection", e)
			}
		} else if !validHost(target) {
			bad("egress %q: use a host name or host:port, without a scheme or path", e)
		}
	}
	// section checks one section of a tab, or of a row's detail.
	var section func(w string, v View, inDetail bool)
	section = func(w string, v View, inDetail bool) {
		m.viewProblems5(w, v, handler, bad)
		if v.Type != "chart" && (v.Chart != "" || v.X != "" || len(v.Series) > 0 || v.Unit != "") {
			bad("%s: chart, x, series and unit are for chart sections", w)
		}
		if v.Detail != nil && v.Type != "table" {
			bad("%s: detail is for tables", w)
		}
		switch v.Type {
		case "table":
			handler(w, v.Source, "read")
			m.wideTableProblems(w, v, bad)
			if len(v.Columns) == 0 {
				bad("%s: a table needs columns", w)
			}
			columns(w, v.Columns, bad)
			fields(w+" filter", v.Filters)
			for i, a := range append(append([]Action{}, v.Toolbar...), v.Actions...) {
				aw := w + " action " + strconv.Quote(a.Label)
				if strings.TrimSpace(a.Label) == "" {
					bad("%s: label is required", aw)
				}
				if h, ok := m.Handlers[a.Handler]; ok && h.Mode == "read" && m.API >= 4 {
					// API 4: a read action opens or downloads, such as an
					// invoice PDF; it changes nothing.
				} else {
					handler(aw, a.Handler, "write")
				}
				af := fields(aw, a.Fields)
				m.actionProblems5(aw, a, i >= len(v.Toolbar), af, bad)
			}
			if v.Detail != nil {
				m.detailProblems(w, v, inDetail, func(dw string, dv View) { section(dw, dv, true) }, bad)
			}
		case "facts":
			handler(w, v.Source, "read")
			if len(v.Items) == 0 {
				bad("%s: facts need items", w)
			}
			columns(w, v.Items, bad)
		case "form":
			handler(w, v.Handler, "")
			if len(v.Fields) == 0 {
				bad("%s: a form needs fields", w)
			}
			fields(w, v.Fields)
		case "view":
			handler(w, v.Source, "read")
			if m.API < 3 {
				bad("%s: view sections need api 3", w)
			}
		case "chart":
			handler(w, v.Source, "read")
			fields(w+" filter", v.Filters)
			m.chartProblems(w, v, bad)
		case "console":
			if _, ok := m.ConsoleOf(v.Console); !ok || m.API < 12 {
				bad("%s: a console section names a declared console (api 12)", w)
			}
		case "frame":
			handler(w, v.Source, "read")
		case "quiet":
			if m.QuietTimes() == "" {
				bad("%s: a quiet section needs contributes.quietTimes", w)
			}
		default:
			bad("%s: type must be table, facts, form, view, chart, console, frame or quiet", w)
		}
	}
	if m.Page != nil {
		text("page title", m.Page.Title, 40)
		if len(m.Page.Tabs) == 0 || len(m.Page.Tabs) > 20 {
			bad("page: declare 1-20 tabs")
		}
		if m.Page.Capabilities != "" {
			handler("page capabilities", m.Page.Capabilities, "read")
			if m.API < 5 {
				bad("page: capabilities need api 5")
			}
		}
		tabs := map[string]bool{}
		for _, t := range m.Page.Tabs {
			where := "tab " + strconv.Quote(t.ID)
			if !tabPattern.MatchString(t.ID) || tabs[t.ID] {
				bad("%s: ids are unique lowercase letters, digits and hyphens", where)
			}
			tabs[t.ID] = true
			if strings.TrimSpace(t.Label) == "" {
				bad("%s: label is required", where)
			}
			if len(t.Sections) == 0 {
				bad("%s: add at least one section", where)
			}
			m.requiresProblems(where, t.Requires, bad)
			for i, v := range t.Sections {
				section(fmt.Sprintf("%s section %d", where, i+1), v, false)
			}
		}
	}
	m.extensionProblems(conn, handler, fields, bad)
	m.api4Problems(handler, fields, bad)
	m.api6Problems(conn, handler, fields, bad)
	m.api15Problems(conn, bad)
	m.api7Problems(files, handler, fields, bad)
	m.api8Problems(files, handler, bad)
	m.areaProblems(bad)
	m.api14Problems(handler, bad)
	m.api10Problems(conn, bad)
	m.api11Problems(conn, bad)
	m.api12Problems(conn, bad)
	if m.Contributes != nil && m.Contributes.WorkIssuePanel != nil && m.API < 13 {
		bad("contributes.workIssuePanel needs api 13")
	}
	m.api16Problems(handler, fields, bad)
	m.api17Problems(files, bad)
	m.api18Problems(bad)
	m.api23Problems(handler, bad)
	m.siteRouteProblems(handler, bad)
	m.signOnProblems(handler, bad)
	m.workCustomerProblems(handler, bad)
	m.networkProblems(handler, bad)
	m.folderProblems(conn, bad)
	m.toolProblems(handler, fields, bad)
	m.searchProblems17(bad)
	m.tourProblems(bad)
	m.tenancyProblems(conn, bad)
	m.layoutProblems(bad)
	m.api25Problems(conn, bad)
	m.api26Problems(handler, bad)
	m.api27Problems(bad)
	m.api28Problems(bad)
	sort.Strings(out)
	return out
}

func columns(where string, list []Column, bad func(string, ...any)) {
	for _, c := range list {
		if c.Key == "" || strings.TrimSpace(c.Label) == "" {
			bad("%s: every column needs a key and a label", where)
		}
		if !formats[c.Format] {
			bad("%s column %q: format must be text, mono, number, bytes, date, status, bool, list, link or meter", where, c.Key)
		}
		for _, t := range c.Tones {
			if !tones[t] {
				bad("%s column %q: tones are good, warn, bad or neutral", where, c.Key)
			}
		}
	}
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func validFile(name string) bool {
	if name == "" || strings.Contains(name, "\\") || path.IsAbs(name) || path.Clean(name) != name || strings.HasPrefix(name, "..") {
		return false
	}
	return strings.HasSuffix(name, ".ts") || strings.HasSuffix(name, ".js")
}

// WildcardHost says whether h is a *.domain egress entry: a domain of at
// least two labels after "*.", with no port.
func WildcardHost(h string) bool {
	d, ok := strings.CutPrefix(h, "*.")
	return ok && strings.Contains(d, ".") && !strings.Contains(d, ":") && validHost(d)
}

// HostMatches says whether host is pattern, or under it when pattern is
// *.domain (at any depth, as credentials' allowed hosts are).
func HostMatches(pattern, host string) bool {
	pattern, host = strings.ToLower(pattern), strings.ToLower(host)
	if d, ok := strings.CutPrefix(pattern, "*."); ok {
		return strings.HasSuffix(host, "."+d)
	}
	return pattern == host
}

func validHost(h string) bool {
	if !hostPattern.MatchString(h) {
		return false
	}
	if host, port, err := net.SplitHostPort(h); err == nil {
		n, _ := strconv.Atoi(port)
		return host != "" && n > 0 && n < 65536
	}
	return true
}

// Validate reports the manifest's problems as one error.
func (m *Manifest) Validate(files map[string]bool) error {
	if p := m.Problems(files); len(p) > 0 {
		return errors.New(strings.Join(p, "; "))
	}
	return nil
}

// Parse reads a manifest, refusing unknown fields so typos are caught.
func Parse(b []byte) (*Manifest, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	var m Manifest
	if err := d.Decode(&m); err != nil {
		return nil, fmt.Errorf("plugin.json: %w", err)
	}
	return &m, nil
}

// Digest is the SHA-256 of the manifest's canonical JSON: what an
// administrator reviewed, compared again when the bundle is installed.
func (m *Manifest) Digest() string {
	b, _ := json.Marshal(m)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// Routes resolves Egress against connection values: the hosts handlers may
// reach and, for each, the environment whose agent relays it. A {field}
// that is empty or not a URL is left out; a via field left empty means the
// host is reached directly.
func (m *Manifest) Routes(values map[string]string) []Route {
	out := []Route{}
	seen := map[string]bool{}
	add := func(r Route) {
		// A host listed twice (two list items) keeps its first route.
		if !seen[strings.ToLower(r.Host)] {
			seen[strings.ToLower(r.Host)] = true
			out = append(out, r)
		}
	}
	for _, e := range m.Egress {
		if rs, ok := m.routes6(e, values); ok {
			for _, r := range rs {
				add(r)
			}
			continue
		}
		target, via, _ := strings.Cut(e, " via ")
		target, pin, _ := strings.Cut(target, " pin ")
		host := target
		if strings.HasPrefix(target, "{") {
			host = URLHost(values[strings.Trim(target, "{}")])
		}
		if host == "" {
			continue
		}
		r := Route{Host: host}
		if via != "" {
			r.Via = strings.TrimSpace(values[strings.Trim(via, "{}")])
		}
		if pin != "" {
			// An empty fingerprint leaves the host to the usual roots.
			r.Pin = Fingerprint(values[strings.Trim(pin, "{}")])
		}
		add(r)
	}
	return out
}

// Hosts lists the hosts of Routes.
func (m *Manifest) Hosts(values map[string]string) []string {
	out := []string{}
	for _, r := range m.Routes(values) {
		out = append(out, r.Host)
	}
	return out
}

// Operations lists the WeManageIt operations the plugin may call.
func (m *Manifest) Operations() []string {
	if m.Permissions == nil {
		return nil
	}
	return m.Permissions.Operations
}

// Writes counts the write handlers.
func (m *Manifest) Writes() int {
	n := 0
	for _, h := range m.Handlers {
		if h.Mode == "write" {
			n++
		}
	}
	return n
}

// CompareVersions orders major.minor.patch versions: -1, 0 or 1.
func CompareVersions(a, b string) int {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < 3; i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}
