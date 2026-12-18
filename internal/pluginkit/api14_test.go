package pluginkit

import (
	"strings"
	"testing"
)

func api14Manifest() Manifest {
	m := api12Manifest()
	m.API = 14
	m.Rights = append(m.Rights, PluginRight{ID: "publish", Label: "Publish apps"})
	m.Handlers["publishOptions"] = Handler{File: "h.ts", Export: "publishOptions", Mode: "read"}
	m.Handlers["publishApply"] = Handler{File: "h.ts", Export: "publishApply", Mode: "write"}
	m.Handlers["publishRemove"] = Handler{File: "h.ts", Export: "publishRemove", Mode: "write"}
	m.Handlers["publishStatus"] = Handler{File: "h.ts", Export: "publishStatus", Mode: "read"}
	m.Handlers["mesh"] = Handler{File: "h.ts", Export: "mesh", Mode: "read"}
	if m.Contributes == nil {
		m.Contributes = &Contributes{}
	}
	m.Contributes.Publish = &Publish{Label: "Reverse proxy", Right: "publish", Options: "publishOptions", Apply: "publishApply", Remove: "publishRemove", Status: "publishStatus"}
	m.Contributes.Mesh = &Mesh{Source: "mesh"}
	return m
}

func TestAPI14Problems(t *testing.T) {
	files := map[string]bool{"h.ts": true}
	good := api14Manifest()
	if p := good.Problems(files); len(p) != 0 {
		t.Fatalf("the example must be valid: %v", p)
	}
	for want, change := range map[string]func(m *Manifest){
		"need api 14":                  func(m *Manifest) { m.API = 13 },
		"publish remove":               func(m *Manifest) { m.Contributes.Publish.Remove = "" },
		"label is required":            func(m *Manifest) { m.Contributes.Publish.Label = "" },
		"which a person needs":         func(m *Manifest) { m.Contributes.Publish.Right = "nope" },
		"publish apply":                func(m *Manifest) { m.Contributes.Publish.Apply = "publishOptions" },
		"contributes.mesh":             func(m *Manifest) { m.Contributes.Mesh.Source = "nope" },
		"without a person to hold":     func(m *Manifest) { h := m.Handlers["publishApply"]; h.Right = "publish"; m.Handlers["publishApply"] = h },
		"runs without a person to ask": func(m *Manifest) { h := m.Handlers["publishApply"]; h.StepUp = true; m.Handlers["publishApply"] = h },
	} {
		m := api14Manifest()
		change(&m)
		p := m.Problems(files)
		if !strings.Contains(strings.Join(p, "\n"), want) {
			t.Errorf("want a problem containing %q, got %v", want, p)
		}
	}
}

// TestCoreContribution: every publish and mesh handler is Core's alone
// (review PX7 1); other handlers and older APIs are not.
func TestCoreContribution(t *testing.T) {
	m := api14Manifest()
	for h, want := range map[string]string{"publishOptions": "publish", "publishApply": "publish", "publishRemove": "publish", "publishStatus": "publish", "mesh": "mesh", "other": "", "": ""} {
		if got := m.CoreContribution(h); got != want {
			t.Errorf("%s: %q, want %q", h, got, want)
		}
	}
	m.API = 13
	if m.CoreContribution("publishApply") != "" {
		t.Error("api 13 has no publish contribution")
	}
}