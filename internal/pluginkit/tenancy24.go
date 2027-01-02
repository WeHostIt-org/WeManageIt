package pluginkit

import (
	"slices"
	"strconv"
)

// Tenancy (plugin API 24) says how the tenants of a WeManageIt use the
// plugin (docs/PLUGINS.md, "Plugins inside tenants"). Without it the plugin
// is the platform's only, whatever an administrator chooses.
//
//   - instanced: each tenant keeps connections of its own, with its own
//     addresses and secrets, and its own storage.
//   - scoped: the platform's connection serves several tenants. An
//     administrator gives each scope (connection.scopes) to at most one of
//     them, and every call for a tenant names one of its scopes.
//
// Only handlers with a tenantRole can be reached from a tenant.
type Tenancy struct {
	Mode string `json:"mode"`
}

// The tenancy modes a manifest may name; a plugin that names none is
// platform only.
const (
	TenantInstanced = "instanced"
	TenantScoped    = "scoped"
)

// TenantRoles are the least tenant roles a handler may ask for.
var TenantRoles = []string{"viewer", "operator", "admin"}

// TenantMode is how tenants use the plugin, "" when they cannot.
func (m *Manifest) TenantMode() string {
	if m.API < 24 || m.Tenancy == nil {
		return ""
	}
	return m.Tenancy.Mode
}

// TenantAllows says whether somebody with role in a tenant may call a
// handler there.
func (m *Manifest) TenantAllows(handler, role string) bool {
	h, ok := m.Handlers[handler]
	need, have := slices.Index(TenantRoles, h.TenantRole), slices.Index(TenantRoles, role)
	return ok && m.TenantMode() != "" && need >= 0 && have >= need
}

// TenantWatches says whether somebody with role in a tenant may watch a
// console there.
func (m *Manifest) TenantWatches(c Console, role string) bool {
	need, have := slices.Index(TenantRoles, c.TenantRole), slices.Index(TenantRoles, role)
	return m.TenantMode() == TenantScoped && need >= 0 && have >= need
}

// platformFieldTypes are connection fields that name something of the
// platform's: its servers, its Shared Values.
var platformFieldTypes = map[string]bool{"agent": true, "sharedValue": true}

func (m *Manifest) tenancyProblems(conn map[string]Field, bad func(string, ...any)) {
	mode := m.TenantMode()
	if m.Tenancy != nil && m.API < 24 {
		bad("tenancy needs api 24")
		return
	}
	switch {
	case m.Tenancy == nil:
	case mode == TenantInstanced:
		if !m.Connection.Multiple {
			bad("tenancy: an instanced plugin keeps several connections (multiple)")
		}
		for id, f := range conn {
			if platformFieldTypes[f.Type] {
				bad("tenancy: connection field %q names something of the platform's (%s), which an instanced plugin's tenants cannot", id, f.Type)
			}
			if len(f.Guards) > 0 {
				bad("tenancy: connection field %q guards handlers, which an instanced plugin's fields cannot", id)
			}
		}
		if len(m.Connection.Folders) > 0 {
			bad("tenancy: an instanced plugin has no connection folders")
		}
	case mode == TenantScoped:
		if m.Connection.Scopes == nil {
			bad("tenancy: a scoped plugin needs connection.scopes")
		}
	default:
		bad("tenancy: mode is instanced or scoped")
	}
	reach := false
	alone := m.ContributionHandlers()
	for name, h := range m.Handlers {
		if h.TenantRole == "" {
			continue
		}
		w := "handler " + strconv.Quote(name)
		reach = true
		switch {
		case m.Tenancy == nil:
			bad("%s: tenantRole needs tenancy", w)
		case !slices.Contains(TenantRoles, h.TenantRole):
			bad("%s: tenantRole is viewer, operator or admin", w)
		case h.Mode != "read" && h.Mode != "write":
			bad("%s: tenantRole is for read and write handlers", w)
		case h.Mode == "write" && h.TenantRole == "viewer":
			bad("%s: a write handler's tenantRole is operator or admin", w)
		case h.Approval != nil || h.NeedsPerson() || h.CallerEmail || h.Bulk != nil:
			bad("%s: a handler with an approval, a right, a switch, a bulk cap, the Change Calendar or callerEmail cannot have a tenantRole", w)
		case alone[name] || m.IsConsoleOpen(name):
			bad("%s: only WeManageIt runs it, so it cannot have a tenantRole", w)
		}
	}
	for _, c := range m.Consoles {
		switch {
		case c.TenantRole == "":
		case mode != TenantScoped:
			bad("console %q: tenantRole needs a scoped plugin", c.ID)
		case !slices.Contains(TenantRoles, c.TenantRole):
			bad("console %q: tenantRole is viewer, operator or admin", c.ID)
		}
	}
	if m.Tenancy != nil && !reach {
		bad("tenancy: give at least one handler a tenantRole")
	}
}

// tenancyGrants: an update that opens the plugin or another of its handlers
// to tenants asks for consent. The Marketplace lists the same (grants.ts).
func (m *Manifest) tenancyGrants() []string {
	mode := m.TenantMode()
	if mode == "" {
		return nil
	}
	out := []string{"tenants:" + mode}
	for name, h := range m.Handlers {
		if h.TenantRole != "" {
			out = append(out, "tenants:"+name+":"+h.TenantRole)
		}
	}
	for _, c := range m.Consoles {
		if c.TenantRole != "" {
			out = append(out, "tenants:console:"+c.ID+":"+c.TenantRole)
		}
	}
	return out
}

// ForTenant is the manifest as somebody with role in a tenant sees it: the
// connection's fields when they keep it, and of the page what their calls
// could fill. Everything about the platform is left out.
func (m *Manifest) ForTenant(role string) Manifest {
	can := func(h string) bool { return h == "" || m.TenantAllows(h, role) }
	out := Manifest{ID: m.ID, Name: m.Name, Version: m.Version, Publisher: m.Publisher, Summary: m.Summary, Description: m.Description,
		Category: m.Category, License: m.License, Homepage: m.Homepage, API: m.API, Icon: m.Icon, Tenancy: m.Tenancy, Egress: []string{}, Handlers: map[string]Handler{}}
	out.Connection = Connection{Fields: []Field{}, Multiple: true}
	if m.TenantMode() == TenantInstanced && role == "admin" {
		out.Connection.Fields, out.Connection.Test, out.Egress = m.Connection.Fields, m.Connection.Test, m.Egress
	}
	for name, h := range m.Handlers {
		if m.TenantAllows(name, role) {
			out.Handlers[name] = Handler{Mode: h.Mode, Label: h.Label, StepUp: h.StepUp, TenantRole: h.TenantRole}
		}
	}
	for _, c := range m.Consoles {
		if m.TenantWatches(c, role) {
			out.Consoles = append(out.Consoles, Console{ID: c.ID, Label: c.Label, TenantRole: c.TenantRole})
		}
	}
	if m.Page == nil {
		return out
	}
	var sections func(list []View) []View
	sections = func(list []View) []View {
		kept := []View{}
		for _, v := range list {
			// Quiet times are about the platform's Servers.
			if v.Type == "quiet" {
				continue
			}
			if c, _ := m.ConsoleOf(v.Console); v.Console != "" && !m.TenantWatches(c, role) || !can(v.Source) || !can(v.Handler) || !can(v.Values) {
				continue
			}
			actions := func(list []Action) []Action {
				return slices.DeleteFunc(slices.Clone(list), func(a Action) bool { return !can(a.Handler) })
			}
			v.Toolbar, v.Actions = actions(v.Toolbar), actions(v.Actions)
			if v.Detail != nil {
				d := *v.Detail
				if d.Sections = sections(d.Sections); len(d.Sections) == 0 {
					v.Detail = nil
				} else {
					v.Detail = &d
				}
			}
			kept = append(kept, v)
		}
		return kept
	}
	page := Page{Title: m.Page.Title, Tabs: []Tab{}}
	if m.Page.Capabilities != "" && can(m.Page.Capabilities) {
		page.Capabilities = m.Page.Capabilities
	}
	for _, t := range m.Page.Tabs {
		if t.Sections = sections(t.Sections); len(t.Sections) > 0 {
			page.Tabs = append(page.Tabs, t)
		}
	}
	out.Page = &page
	return out
}
