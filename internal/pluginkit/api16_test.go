package pluginkit

import (
	"encoding/json"
	"testing"
)

// TestWorkExtensions covers the manifest checks of plugin API 16.
func TestWorkExtensions(t *testing.T) {
	load := func(api int, edit func(c *Contributes)) Manifest {
		var m Manifest
		_ = json.Unmarshal([]byte(extended), &m)
		m.API = api
		m.Contributes.ProcedureSteps, m.Contributes.SyncKinds = nil, nil
		m.Contributes.WorkFieldTypes = []WorkFieldType{{ID: "serial", Label: "Serial", Validate: "overview"}}
		m.Contributes.WorkCardBadges = &WorkCardBadges{Label: "Deploys", Source: "overview"}
		m.Contributes.WorkGadgets = []WorkGadget{{ID: "deploys", Label: "Deploys", Source: "overview"}}
		m.Contributes.WorkRequestForms = []WorkRequestForm{{ID: "access", Label: "Access", Validate: "overview", Fields: []Field{{ID: "team", Label: "Team", Type: "text"}}}}
		if edit != nil {
			edit(m.Contributes)
		}
		return m
	}
	files := map[string]bool{"main.ts": true}
	if m := load(16, nil); len(m.Problems(files)) != 0 {
		t.Fatalf("valid extensions: %v", m.Problems(files))
	}
	bad := map[string]Manifest{
		"api 15":         load(15, nil),
		"write handler":  load(16, func(c *Contributes) { c.WorkGadgets[0].Source = "release" }),
		"no handler":     load(16, func(c *Contributes) { c.WorkFieldTypes[0].Validate = "nope" }),
		"duplicate id":   load(16, func(c *Contributes) { c.WorkGadgets = append(c.WorkGadgets, c.WorkGadgets[0]) }),
		"bad id":         load(16, func(c *Contributes) { c.WorkFieldTypes[0].ID = "Not Valid" }),
		"long label":     load(16, func(c *Contributes) { c.WorkCardBadges.Label = "A label that is far too long for a card badge source" }),
		"no form fields": load(16, func(c *Contributes) { c.WorkRequestForms[0].Fields = nil }),
		"secret field": load(16, func(c *Contributes) {
			c.WorkRequestForms[0].Fields = []Field{{ID: "pw", Label: "Password", Type: "secret"}}
		}),
		"options handler": load(16, func(c *Contributes) {
			c.WorkRequestForms[0].Fields = []Field{{ID: "team", Label: "Team", Type: "select", OptionsFrom: "overview"}}
		}),
		"write validator": load(16, func(c *Contributes) { c.WorkRequestForms[0].Validate = "release" }),
	}
	for name, m := range bad {
		if p := m.Problems(files); len(p) == 0 {
			t.Errorf("%s: expected a problem", name)
		}
	}
}
