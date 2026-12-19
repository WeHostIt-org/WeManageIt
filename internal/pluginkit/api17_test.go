package pluginkit

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// TestFlowTemplatesManifest: an API 17 plugin lists its Flow templates by
// ID and file; each file must be a .json file of the bundle, IDs are
// unique, an older API may not list them, and each template is named in
// the plugin's grants so an update that adds one is reviewed.
func TestFlowTemplatesManifest(t *testing.T) {
	m := Manifest{ID: "dev.example.panel", Name: "Panel", Version: "1.0.0", API: 17, Summary: "A panel.",
		Contributes: &Contributes{FlowTemplates: []FlowTemplateRef{{ID: "safe-restart", File: "templates/safe-restart.json"}}}}
	var bad []string
	add := func(f string, a ...any) { bad = append(bad, f) }
	m.api17Problems(map[string]bool{"templates/safe-restart.json": true}, add)
	if len(bad) != 0 {
		t.Fatalf("a valid template: %v", bad)
	}
	if g := m.grants17(); !slices.Equal(g, []string{"flow-template:safe-restart"}) {
		t.Fatalf("grants %v", g)
	}
	for name, c := range map[string]struct {
		api  int
		list []FlowTemplateRef
		want string
	}{
		"older api":    {16, []FlowTemplateRef{{ID: "a", File: "a.json"}}, "needs api 17"},
		"bad id":       {17, []FlowTemplateRef{{ID: "Bad ID", File: "a.json"}}, "id is lowercase"},
		"twice":        {17, []FlowTemplateRef{{ID: "a", File: "a.json"}, {ID: "a", File: "a.json"}}, "listed twice"},
		"not json":     {17, []FlowTemplateRef{{ID: "a", File: "a.ts"}}, ".json file"},
		"outside":      {17, []FlowTemplateRef{{ID: "a", File: "../a.json"}}, ".json file"},
		"not in there": {17, []FlowTemplateRef{{ID: "a", File: "b.json"}}, "is not in the bundle"},
	} {
		bad = nil
		m.API, m.Contributes.FlowTemplates = c.api, c.list
		m.api17Problems(map[string]bool{"a.json": true}, add)
		if !slices.ContainsFunc(bad, func(s string) bool { return strings.Contains(s, c.want) }) {
			t.Errorf("%s: %v, want %q", name, bad, c.want)
		}
	}
}

const formLoginManifest = `{"id":"dev.example.vault","name":"Vault","version":"1.0.0","publisher":"Example","summary":"API 17 fixture","category":"other","license":"MIT","api":17,
 "connection":{"multiple":true,"fields":[{"id":"url","label":"Address","type":"url","required":true},
   {"id":"user","label":"User","type":"text"},{"id":"token","label":"Admin Token","type":"secret","required":true}],
  "auth":[{"host":"{url}","type":"form-login","ttl":"20m","form":{"url":"{url}/admin","body":{"token":"{token}","user":"{user}"},"cookies":["VW_ADMIN"]}}]},
 "egress":["{url}"],
 "handlers":{"list":{"file":"main.ts","export":"list","mode":"read"}},
 "page":{"title":"Vault","tabs":[{"id":"users","label":"Users","sections":[{"type":"table","title":"Users","source":"list","connections":"all","columns":[{"key":"email","label":"Email"}]}]}]},
 "contributes":{"search":[{"type":"user","label":"Users","mode":"live","handler":"list","perConnection":true}]}}`

// TestAPI17Manifest: a form-login credential sends its form to its own
// host, names a secret and the cookies it keeps; a table may read every
// connection and a live search type run per connection, only for plugins
// with several connections; host backups.read needs API 17.
func TestAPI17Manifest(t *testing.T) {
	files := map[string]bool{"main.ts": true}
	load := func(edit func(m *Manifest)) Manifest {
		var m Manifest
		if err := json.Unmarshal([]byte(formLoginManifest), &m); err != nil {
			t.Fatal(err)
		}
		if edit != nil {
			edit(&m)
		}
		return m
	}
	if v := load(nil); len(v.Problems(files)) != 0 {
		t.Fatalf("valid: %v", v.Problems(files))
	}
	v := load(nil)
	if held := v.HeldFields(); !held["token"] || !held["user"] || held["url"] {
		t.Fatalf("held fields %v", held)
	}
	for name, c := range map[string]struct {
		edit func(m *Manifest)
		want string
	}{
		"older api":     {func(m *Manifest) { m.API = 16 }, "form-login needs api 17"},
		"no form":       {func(m *Manifest) { m.Connection.Auth[0].Form = nil }, "form-login needs form"},
		"other host":    {func(m *Manifest) { m.Connection.Auth[0].Form.URL = "https://evil.example/admin" }, "the entry's host followed by a path"},
		"dot segments":  {func(m *Manifest) { m.Connection.Auth[0].Form.URL = "{url}/../admin" }, "the entry's host followed by a path"},
		"no secret":     {func(m *Manifest) { m.Connection.Auth[0].Form.Body = map[string]string{"user": "{user}"} }, "at least one secret"},
		"unknown field": {func(m *Manifest) { m.Connection.Auth[0].Form.Body["x"] = "{nope}" }, "not a connection field"},
		"no cookies":    {func(m *Manifest) { m.Connection.Auth[0].Form.Cookies = nil }, "1 to 10 cookies"},
		"bad cookie":    {func(m *Manifest) { m.Connection.Auth[0].Form.Cookies = []string{"a b"} }, "not a cookie name"},
		"bad method":    {func(m *Manifest) { m.Connection.Auth[0].Form.Method = "GET" }, "POST or PUT"}, "empty success": {func(m *Manifest) { m.Connection.Auth[0].Form.Success = &FormSuccess{} }, "names a status or a cookie"},
		"success 401":    {func(m *Manifest) { m.Connection.Auth[0].Form.Success = &FormSuccess{Status: []int{401}} }, "not a 2xx or 3xx"},
		"success cookie": {func(m *Manifest) { m.Connection.Auth[0].Form.Success = &FormSuccess{Cookie: "other"} }, "not one of the form's cookies"},
		"form elsewhere": {func(m *Manifest) { m.Connection.Auth[0].Type, m.Connection.Auth[0].Token = "bearer", "{token}" }, "form is for form-login"},
		"path":           {func(m *Manifest) { m.Connection.Auth[0].Path = "/admin/" }, "takes no path"},
		"one connection": {func(m *Manifest) { m.Connection.Multiple = false }, "plugins with several connections"},
		"paged":          {func(m *Manifest) { m.Page.Tabs[0].Sections[0].Paging = "server" }, "is not paged"},
		"other value":    {func(m *Manifest) { m.Page.Tabs[0].Sections[0].Connections = "some" }, "connections is all"},
		"indexed search": {func(m *Manifest) { m.Contributes.Search[0].Mode = "" }, "perConnection is for live types"},
		"backups api 16": {func(m *Manifest) { m.API, m.Host = 16, []string{"backups.read"} }, "backups.read needs api 17"},
	} {
		v := load(c.edit)
		p := v.Problems(files)
		if !slices.ContainsFunc(p, func(s string) bool { return strings.Contains(s, c.want) }) {
			t.Errorf("%s: %v, want %q", name, p, c.want)
		}
	}
}
