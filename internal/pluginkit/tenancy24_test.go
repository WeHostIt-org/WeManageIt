package pluginkit

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func tenancyManifest(t *testing.T, change func(m map[string]any)) (*Manifest, string) {
	t.Helper()
	raw := map[string]any{}
	if err := json.Unmarshal([]byte(`{"id":"dev.example.t","name":"T","version":"1.0.0","publisher":"E","summary":"s","category":"cloud","license":"MIT","api":24,
 "tenancy":{"mode":"instanced"},"egress":["{url}"],
 "connection":{"multiple":true,"test":"view","fields":[{"id":"url","label":"Address","type":"url"}]},
 "handlers":{"view":{"file":"h.ts","export":"view","mode":"read","tenantRole":"viewer"},"change":{"file":"h.ts","export":"change","mode":"write","tenantRole":"operator","label":"Change"},"own":{"file":"h.ts","export":"own","mode":"read"}},
 "page":{"title":"T","tabs":[{"id":"a","label":"A","sections":[
  {"type":"facts","title":"F","source":"view","items":[{"key":"k","label":"K"}],"actions":[{"label":"Change","handler":"change"}]},
  {"type":"facts","title":"O","source":"own","items":[{"key":"k","label":"K"}]}]}]}}`), &raw); err != nil {
		t.Fatal(err)
	}
	if change != nil {
		change(raw)
	}
	b, _ := json.Marshal(raw)
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	err := m.Validate(nil)
	if err == nil {
		return &m, ""
	}
	return &m, err.Error()
}

// TestTenancyManifest checks what a manifest may say about tenants, and
// that what it opens to them asks for consent.
func TestTenancyManifest(t *testing.T) {
	m, problem := tenancyManifest(t, nil)
	if problem != "" {
		t.Fatal(problem)
	}
	for _, g := range []string{"tenants:instanced", "tenants:view:viewer", "tenants:change:operator"} {
		if !slices.Contains(m.Grants(), g) {
			t.Errorf("no grant %s in %v", g, m.Grants())
		}
	}
	handler := func(m map[string]any, name string) map[string]any {
		return m["handlers"].(map[string]any)[name].(map[string]any)
	}
	tab := func(m map[string]any) map[string]any {
		return m["page"].(map[string]any)["tabs"].([]any)[0].(map[string]any)
	}
	section := func(m map[string]any) map[string]any { return tab(m)["sections"].([]any)[0].(map[string]any) }
	field := func(f map[string]any) func(map[string]any) {
		return func(m map[string]any) {
			c := m["connection"].(map[string]any)
			c["fields"] = append(c["fields"].([]any), f)
		}
	}
	for want, change := range map[string]func(map[string]any){
		"tenancy needs api 24":                            func(m map[string]any) { m["api"] = 23 },
		"mode is instanced or scoped":                     func(m map[string]any) { m["tenancy"] = map[string]any{"mode": "both"} },
		"tenantRole needs tenancy":                        func(m map[string]any) { delete(m, "tenancy") },
		"needs connection.scopes":                         func(m map[string]any) { m["tenancy"] = map[string]any{"mode": "scoped"} },
		"keeps several connections":                       func(m map[string]any) { m["connection"].(map[string]any)["multiple"] = false },
		"tenantRole is viewer, operator":                  func(m map[string]any) { handler(m, "view")["tenantRole"] = "owner" },
		"write handler's tenantRole":                      func(m map[string]any) { handler(m, "change")["tenantRole"] = "viewer" },
		"for read and write handlers":                     func(m map[string]any) { handler(m, "change")["mode"] = "job" },
		"cannot have a tenantRole":                        func(m map[string]any) { handler(m, "change")["change"] = true },
		"something of the platform's":                     field(map[string]any{"id": "server", "label": "Server", "type": "agent"}),
		"console \"c\": tenantRole needs a scoped plugin": func(m map[string]any) { m["consoles"] = []any{map[string]any{"id": "c", "tenantRole": "viewer"}} },
		"card title names a column":                       func(m map[string]any) { section(m)["card"] = map[string]any{"title": "x"} },
		"card is for tables":                              func(m map[string]any) { section(m)["card"] = map[string]any{"title": "x"} },
		"refresh is 30-3600":                              func(m map[string]any) { section(m)["refresh"] = 5 },
		"sections of a detail page":                       func(m map[string]any) { section(m)["tab"] = "Console" },
		"tenantsOnly needs tenancy":                       func(m map[string]any) { delete(m, "tenancy"); tab(m)["tenantsOnly"] = true },
		"and tenantsOnly need api 24":                     func(m map[string]any) { m["api"] = 23; section(m)["refresh"] = 60 },
		"at least one handler": func(m map[string]any) {
			delete(handler(m, "view"), "tenantRole")
			delete(handler(m, "change"), "tenantRole")
		},
	} {
		if _, problem := tenancyManifest(t, change); !strings.Contains(problem, want) {
			t.Errorf("want a problem with %q, got %q", want, problem)
		}
	}
}

// TestTenancyRoles checks who may call what, and what of the manifest a
// role in a tenant sees.
func TestTenancyRoles(t *testing.T) {
	m, _ := tenancyManifest(t, nil)
	for _, c := range []struct {
		handler, role string
		want          bool
	}{{"view", "viewer", true}, {"view", "admin", true}, {"change", "viewer", false}, {"change", "operator", true}, {"own", "admin", false}, {"none", "admin", false}, {"view", "", false}} {
		if got := m.TenantAllows(c.handler, c.role); got != c.want {
			t.Errorf("%s calls %s: %v", c.role, c.handler, got)
		}
	}
	v, a := m.ForTenant("viewer"), m.ForTenant("admin")
	if len(v.Handlers) != 1 || len(v.Connection.Fields) != 0 || len(v.Egress) != 0 || len(v.Page.Tabs[0].Sections) != 1 || len(v.Page.Tabs[0].Sections[0].Actions) != 0 {
		t.Errorf("a viewer sees %+v", v)
	}
	if len(a.Handlers) != 2 || len(a.Connection.Fields) != 1 || len(a.Page.Tabs[0].Sections) != 1 || len(a.Page.Tabs[0].Sections[0].Actions) != 1 {
		t.Errorf("an admin sees %+v", a)
	}
	if len(m.Page.Tabs[0].Sections) != 2 || len(m.Page.Tabs[0].Sections[0].Actions) != 1 {
		t.Error("trimming for a tenant changed the manifest itself")
	}
	m.Page.Tabs = append(m.Page.Tabs, Tab{ID: "quiet", Label: "Quiet Times", Sections: []View{{Type: "quiet"}}})
	if q := m.ForTenant("admin"); len(q.Page.Tabs) != 1 {
		t.Errorf("a tenant sees the platform's quiet times: %+v", q.Page.Tabs)
	}
	m.API = 23
	if m.TenantAllows("view", "admin") {
		t.Error("an older manifest reaches a tenant")
	}
}
